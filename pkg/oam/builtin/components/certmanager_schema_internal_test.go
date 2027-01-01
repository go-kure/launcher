package components

import (
	"reflect"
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

// withoutSetsAt copies each node on the way to a path and below it: the schema
// it is given keeps its sets.
func TestWithoutSetsAt_LeavesItsInput(t *testing.T) {
	build := func() map[string]oam.PropertySchema {
		leaf := func() *oam.PropertySchema {
			return &oam.PropertySchema{Type: oam.PropertyTypeString, Enum: []any{"a"}}
		}
		template := oam.PropertySchema{Type: oam.PropertyTypeObject, Properties: map[string]oam.PropertySchema{
			"field": *leaf(),
			"list":  {Type: oam.PropertyTypeArray, Items: leaf()},
			"map":   {Type: oam.PropertyTypeObject, AdditionalPropertiesSchema: leaf()},
		}}
		solver := oam.PropertySchema{Type: oam.PropertyTypeObject, Properties: map[string]oam.PropertySchema{"template": template}}
		return map[string]oam.PropertySchema{"solvers": {Type: oam.PropertyTypeArray, Items: &solver}}
	}
	in := build()
	out := withoutSetsAt(in, []string{"solvers[].template"})
	if !reflect.DeepEqual(in, build()) {
		t.Error("withoutSetsAt wrote into the schema it was given")
	}
	got := out["solvers"].Items.Properties["template"].Properties
	if got["field"].Enum != nil || got["list"].Items.Enum != nil || got["map"].AdditionalPropertiesSchema.Enum != nil {
		t.Errorf("a set is left below the path: %+v", got)
	}
}

// launcherRequired are the fields published required that the kind reads
// itself, by path: no CRD says them.
var launcherRequired = map[string][]string{
	"ocirepository": {"url"},
	"helmrelease":   {"endpoints[].port", "endpoints[].selector", "endpoints[].selector.matchLabels"},
}

// Every other field published required below the cert-manager, Flux and
// mariadb-operator job kinds is one their CRD requires: the required lists of the Kubernetes types they hold
// (apiRequired) add none the API does not ask for.
func TestSchemas_RequireOnlyWhatTheCRDRequires(t *testing.T) {
	t.Parallel()
	for component, c := range map[string]struct {
		handler oam.PropertySchemaProvider
		// floor is what the walk meets today: a walk that reaches less proves
		// less.
		floor int
	}{
		"certificate":              {&CertificateHandler{}, 2},
		"clusterissuer":            {&ClusterIssuerHandler{}, 2},
		"issuer":                   {&IssuerHandler{}, 2},
		"artifactgenerator":        {&ArtifactGeneratorHandler{}, 9},
		"bucket":                   {&BucketHandler{}, 9},
		"fluxcd-alert":             {&FluxcdAlertHandler{}, 5},
		"fluxcd-kustomization":     {&FluxcdKustomizationHandler{}, 17},
		"fluxcd-provider":          {&FluxcdProviderHandler{}, 4},
		"fluxcd-receiver":          {&FluxcdReceiverHandler{}, 11},
		"gitrepository":            {&GitRepositoryHandler{}, 7},
		"helmchart":                {&HelmChartHandler{}, 7},
		"helmrelease":              {&HelmReleaseHandler{}, 28},
		"helmrepository":           {&HelmRepositoryHandler{}, 4},
		"imagepolicy":              {&ImagePolicyHandler{}, 4},
		"imagerepository":          {&ImageRepositoryHandler{}, 6},
		"imageupdateautomation":    {&ImageUpdateAutomationHandler{}, 12},
		"ocirepository":            {&OCIRepositoryHandler{}, 8},
		"resourcesetinputprovider": {&ResourceSetInputProviderHandler{}, 8},

		"mariadb":                {&MariadbHandler{}, 225},
		"mariadb-backup":         {&MariadbBackupHandler{}, 46},
		"mariadb-physicalbackup": {&MariadbPhysicalBackupHandler{}, 31},
		"mariadb-restore":        {&MariadbRestoreHandler{}, 42},
		"mariadb-sqljob":         {&MariadbSqlJobHandler{}, 27},

		"replicationdestination": {&ReplicationDestinationHandler{}, 142},
		"replicationsource":      {&ReplicationSourceHandler{}, 192},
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
					if !slices.Contains(crd.Required, name) && !slices.Contains(launcherRequired[component], path+name) {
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
		walk("", oam.PropertySchema{Properties: c.handler.PropertySchema()}, spec)
		if required < c.floor {
			t.Errorf("%s: the walk met %d required fields, want %d or more", component, required, c.floor)
		}
	}
}
