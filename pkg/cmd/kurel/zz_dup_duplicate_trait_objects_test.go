package kurel

func duplicateApp(webComponent, shapeComponents, policies string) string {
	return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: default
spec:
  components:
` + webComponent + shapeComponents + policies
}
