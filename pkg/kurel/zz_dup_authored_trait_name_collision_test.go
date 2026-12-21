package kurel

const (
	scalerTrait = `        - type: scaler
          properties:
            minReplicas: 2
            maxReplicas: 4
            enablePDB: true
`
	rbacTrait = `        - type: rbac
          properties:
            clusterWide: true
            rules:
              - apiGroups: [""]
                resources: [pods]
                verbs: [get]
`
	networkPolicyTrait = `        - type: networkpolicy
          properties:
            ingress: []
`
)
