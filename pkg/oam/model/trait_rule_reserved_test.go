package model_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// A trait a `kind: Trait` document emits, on a part or on the carrier, is held
// to the platform-reserved keys (go-kure/launcher#2076). Its parts are not, as
// a Model document's are not.

// routedCarrier is a component that carries the trait and has a service port.
func routedCarrier() []oam.Component {
	return []oam.Component{{
		Name: "web", Type: "webservice",
		Properties: map[string]any{"image": "nginx:1.27", "port": 80},
		Traits:     []oam.Trait{{Type: stampType}},
	}}
}

func TestTraitRule_ReservedKeyOnAnEmittedTraitIsRefused(t *testing.T) {
	const carrier = `  components: []
  carrierTraits:
    - id: route
      type: %TYPE%
      properties:
        %PROPS%
        rules: [%RULE%]
`
	doc := func(typ, props, rule string) string {
		return strings.NewReplacer("%TYPE%", typ, "%PROPS%", props, "%RULE%", rule).Replace(carrier)
	}
	const part = `  components:
    - id: extra
      name: extra
      type: webservice@v1
      properties: {image: "nginx:1.27", port: 80}
      traits:
        - type: httproute.launcher.gokure.dev@v1
          properties:
            platformClass: {name: other, namespace: infra}
            rules: [{}]
`
	for _, tc := range []struct{ name, body, key string }{
		{"carrier platformClass", doc("httproute.launcher.gokure.dev@v1", "platformClass: {name: other, namespace: infra}\n        servicePort: 80", "{}"), "platformClass"},
		{"carrier networkPolicy", doc("ingress.launcher.gokure.dev@v1", "networkPolicy: {trafficSources: []}\n        servicePort: 80", "{host: app.example.com, paths: [{}]}"), "networkPolicy"},
		{"part platformClass", part, "platformClass"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr, _ := registeredTrait(t, traitHeader+tc.body)
			_, err := objects(t, tr, routedCarrier(), nil)
			if err == nil || !strings.Contains(err.Error(), tc.key) || !strings.Contains(err.Error(), "platform-reserved") {
				t.Fatalf("error = %v, want the refusal of %s", err, tc.key)
			}
		})
	}
}

// A part keeps the keys its Component Kind reserves, and `expose` writes its
// own reserved values on the trait it emits.
func TestTraitRule_WhatStaysAllowed(t *testing.T) {
	t.Run("part with nodeSelector", func(t *testing.T) {
		tr, _ := registeredTrait(t, traitHeader+`  components:
    - id: extra
      name: extra
      type: webservice@v1
      properties: {image: "nginx:1.27", port: 80, nodeSelector: {disk: ssd}}
`)
		objectsOK(t, tr, routedCarrier(), nil)
	})
	t.Run("carrier expose", func(t *testing.T) {
		tr, _ := registeredTrait(t, traitHeader+`  components: []
  carrierTraits:
    - id: route
      type: expose.launcher.gokure.dev@v1
      properties: {hostnames: [app.example.com], servicePort: 80}
`)
		app := &oam.Application{
			APIVersion: oam.SupportedAPIVersion, Kind: "Application",
			Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
			Spec:     oam.ApplicationSpec{Components: routedCarrier()},
		}
		ctx := oam.TransformContext{Namespace: "demo", Classes: []oam.ClusterClass{{
			Name: "nginx", Type: "networking.k8s.io/v1/IngressClass", Default: true,
			TrafficFrom: []oam.ClusterTrafficSource{{Namespace: "ingress-nginx"}},
		}}}
		if _, err := tr.Transform(app, ctx); err != nil {
			t.Fatalf("Transform: %v", err)
		}
	})
}
