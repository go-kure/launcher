package components

import (
	"slices"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"

	"github.com/go-kure/launcher/pkg/oam"
)

// The solver's pod template is made of the types a pod is made of, and the two
// issuer kinds share one Go type: taking the sets off their schemas writes into
// no node a pod's schema holds.
func TestCertManagerSchemas_DroppedSetsStayOnPods(t *testing.T) {
	(&IssuerHandler{}).schema()
	(&ClusterIssuerHandler{}).schema()

	tolerations := (&DeploymentHandler{}).schema()["template"].Properties["spec"].Properties["tolerations"]
	if tolerations.Items == nil || len(tolerations.Items.Properties["operator"].Enum) == 0 {
		t.Errorf("deployment template.spec.tolerations[].operator publishes no set: %+v", tolerations)
	}
}

// Every field published required below the cert-manager kinds is one their CRD
// requires, so the required lists of the Kubernetes types a solver's pod
// template holds (apiRequired) add none the API does not ask for.
func TestCertManagerSchemas_RequireOnlyWhatTheCRDRequires(t *testing.T) {
	for component, h := range map[string]oam.PropertySchemaProvider{
		"certificate":   &CertificateHandler{},
		"clusterissuer": &ClusterIssuerHandler{},
		"issuer":        &IssuerHandler{},
	} {
		var spec apiextensionsv1.JSONSchemaProps
		for _, version := range generatedKindCRDOf(t, component).Spec.Versions {
			if version.Name == generatedKindCRDVersion(component) {
				spec = version.Schema.OpenAPIV3Schema.Properties["spec"]
			}
		}
		required := 0
		var walk func(path string, node oam.PropertySchema, crd apiextensionsv1.JSONSchemaProps)
		walk = func(path string, node oam.PropertySchema, crd apiextensionsv1.JSONSchemaProps) {
			for name, field := range node.Properties {
				child := crd.Properties[name]
				if field.Required {
					required++
					if !slices.Contains(crd.Required, name) {
						t.Errorf("%s: %s%s is published required, and its CRD does not require it", component, path, name)
					}
				}
				if field.Items != nil {
					var items apiextensionsv1.JSONSchemaProps
					if child.Items != nil && child.Items.Schema != nil {
						items = *child.Items.Schema
					}
					walk(path+name+"[].", *field.Items, items)
					continue
				}
				walk(path+name+".", field, child)
			}
		}
		walk("", oam.PropertySchema{Properties: h.PropertySchema()}, spec)
		// A walk that reaches nothing proves nothing.
		if required < 2 {
			t.Errorf("%s: the walk met %d required fields", component, required)
		}
	}
}
