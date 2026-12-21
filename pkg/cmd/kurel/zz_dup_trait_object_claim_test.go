package kurel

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
