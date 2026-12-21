package kurel

// postgresqlRecoveryApp is a postgresql component recovered from an inline
// object store, so that it emits the recovery ObjectStore beside its Cluster,
// with a pooler, followed by traitsYAML (indented for the component's traits
// list), and a webservice, then extraComponentsYAML (more components, or
// empty) and policiesYAML (for spec.policies, or empty).
func postgresqlRecoveryApp(traitsYAML, extraComponentsYAML, policiesYAML string) string {
	return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: shop
spec:
  components:
    - name: db
      type: postgresql
      properties:
        pooler:
          enabled: true
        recovery:
          source:
            serverName: origin
            objectStore:
              destinationPath: s3://bucket/origin/
              s3Credentials:
                inheritFromIAMRole: true
      traits:
` + traitsYAML + `    - name: api
      type: webservice
      properties:
        image: ghcr.io/example/api:v1.0.0
        port: 9090
` + extraComponentsYAML + policiesYAML
}
