package kurel

// helmNamesApp is a document named shop, in namespace default, holding
// components.
func helmNamesApp(components string) string {
	return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: default
spec:
  components:
` + components
}
