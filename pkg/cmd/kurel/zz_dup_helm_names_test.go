package kurel

import (
	helmv2 "github.com/fluxcd/helm-controller/api/v2"
)

// The defaults of namingChart's three names. Each ends in the digest of what it
// names, so these also pin that a change of go-kure/launcher#787 moved none.
// The values ConfigMap and Secret end in the first ten hex digits of the sha256
// of their stored YAML ("replicaCount: 2\n" and "password: not-a-real-one\n");
// go-kure/launcher#1639 moved them when the bytes changed from JSON to YAML.
const (
	chartSourceDefault    = "shop-source-d3f34901c4"
	chartConfigMapDefault = "chart-values-e15c415d62"
	chartSecretDefault    = "chart-secret-values-4771132499"
)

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

// namingChart is a helm component with an inline source, a values ConfigMap and
// a values Secret: the names the helm rule resolves.
const namingChart = `    - name: chart
      type: helm
      properties:
        chart: podinfo
        source:
          url: https://charts.example.com
        valuesMode: configMap
        values:
          replicaCount: 2
        secretValues:
          password: not-a-real-one
`

// releaseNames lists what hr reads by name: its chart source, then each
// valuesFrom entry, as "Kind/name".
func releaseNames(hr *helmv2.HelmRelease) []string {
	var out []string
	if hr.Spec.Chart != nil {
		out = append(out, hr.Spec.Chart.Spec.SourceRef.Kind+"/"+hr.Spec.Chart.Spec.SourceRef.Name)
	}
	if hr.Spec.ChartRef != nil {
		out = append(out, hr.Spec.ChartRef.Kind+"/"+hr.Spec.ChartRef.Name)
	}
	for _, from := range hr.Spec.ValuesFrom {
		out = append(out, from.Kind+"/"+from.Name)
	}
	return out
}
