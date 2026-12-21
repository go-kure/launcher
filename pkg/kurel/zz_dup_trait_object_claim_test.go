package kurel

import (
	"testing"
)

// buildErr builds components with the test cluster profile and returns the
// build's own verdict.
func buildErr(t *testing.T, components string) error {
	t.Helper()
	_, err := buildWithProfile(t, duplicateApp(components, "", ""), testClusterYAML)
	return err
}

// claimCiliumTrait is a cilium-networkpolicy trait, whose `name` is required.
func claimCiliumTrait(name string) string {
	return `        - type: cilium-networkpolicy
          properties:
            name: ` + name + `
            endpointSelector: {}
            ingress:
              - fromEndpoints:
                  - matchLabels:
                      app: frontend
`
}

const (
	claimIngressTrait = `        - type: ingress
          properties:
            rules:
              - host: shop.example.com
                paths:
                  - path: /
`
	claimHTTPRouteTrait = `        - type: httproute
          properties:
            parentRefs:
              - name: gw
            rules:
              - backendRefs:
                  - port: 8080
`
	// claimVolSyncTrait backs up claim "data": its ReplicationSource's default
	// name is "data-backup", whichever component carries it.
	claimVolSyncTrait = `        - type: volsync
          properties:
            sourcePVC: data
            schedule: "0 2 * * *"
`
	// claimMonitoringTrait scrapes the component's Service: its VMServiceScrape's
	// default name is the component's own.
	claimMonitoringTrait = `        - type: monitoring
          properties:
            interval: 30s
`
)

// claimWorkload is a webservice component carrying traits.
func claimWorkload(name, traits string) string {
	return `    - name: ` + name + `
      type: webservice
      properties:
        image: ghcr.io/example/` + name + `:v1.0.0
        port: 8080
      traits:
` + traits
}
