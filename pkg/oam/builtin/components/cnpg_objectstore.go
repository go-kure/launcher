package components

import (
	barmanv1 "github.com/cloudnative-pg/plugin-barman-cloud/api/v1"
	kurecnpg "github.com/go-kure/kure/pkg/kubernetes/cnpg"
	"github.com/go-kure/kure/pkg/stack"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// CnpgObjectStoreHandler handles OAM cnpg-objectstore components: the
// kind-named, full-fidelity projection of a Barman Cloud plugin
// barmancloud.cnpg.io/v1 ObjectStore, the backup and WAL archive destination a
// CloudNativePG Cluster references through the plugin.
//
// Its properties are exactly the top-level fields of barmanv1.ObjectStoreSpec,
// under their json names, decoded strictly as cnpg-cluster's are, and the
// handler adds nothing to what was authored: unlike postgresql's object store
// it derives no credential key names of its own.
// TestCnpgObjectStoreSchema_CoversObjectStoreSpec keeps the published key set
// equal to the upstream json tags.
type CnpgObjectStoreHandler struct{}

// CanHandle returns true for the cnpg-objectstore component type.
func (h *CnpgObjectStoreHandler) CanHandle(componentType string) bool {
	return componentType == "cnpg-objectstore"
}

// PropertySchema declares every top-level barmanv1.ObjectStoreSpec field by
// its json name, with the fields of each below it (withAPIDepth), less the
// server name the kind refuses.
func (h *CnpgObjectStoreHandler) PropertySchema() map[string]oam.PropertySchema {
	return derivedSchema("cnpg-objectstore", h.schema)
}

// schema derives what PropertySchema publishes.
func (h *CnpgObjectStoreHandler) schema() map[string]oam.PropertySchema {
	return withAPIDepth("cnpg-objectstore", publishNestedRequired("cnpg-objectstore", h.declaredSchema()))
}

// declaredSchema is PropertySchema before publishNestedRequired.
func (h *CnpgObjectStoreHandler) declaredSchema() map[string]oam.PropertySchema {
	const ref = " Decoded strictly into the Barman Cloud plugin API type: see the ObjectStoreSpec reference in the plugin's documentation for its fields."
	return oam.DeclareBounds(map[string]oam.PropertySchema{
		"configuration":                {Type: oam.PropertyTypeObject, AdditionalProperties: true, Required: true, Description: "Required. The object store: destinationPath (required), endpointURL, the s3Credentials, azureCredentials or googleCredentials, and the wal and data backup settings." + ref},
		"retentionPolicy":              {Type: oam.PropertyTypeString, Description: "How long backups are kept, as <n><d|w|m> (for example 30d)."},
		"instanceSidecarConfiguration": {Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: "Configuration of the plugin sidecar in the Cluster's instance pods: env, resources, retentionPolicyIntervalSeconds, additionalContainerArgs, logLevel. A policy cpu/memory maximum caps its resources." + ref},
	}, cnpgObjectStoreBounds())
}

// cnpgObjectStoreDefaultedZeroFields lists the ObjectStoreSpec fields on which
// an authored 0, false or "" would be silently replaced, keyed and valued as
// cnpgClusterDefaultedZeroFields is. TestCnpgKindsDefaultedZeroFields_MatchCRD
// derives it from the linked Barman Cloud plugin module.
var cnpgObjectStoreDefaultedZeroFields = map[string]string{
	"instanceSidecarConfiguration.logLevel":                       `"info"`,
	"instanceSidecarConfiguration.retentionPolicyIntervalSeconds": "1800",
}

// ToApplicationConfig decodes an OAM cnpg-objectstore component into a
// CnpgObjectStoreConfig, under the same null contract and strict decode as
// cnpg-cluster. configuration.destinationPath, which the ObjectStore CRD
// requires, must be authored and non-empty: the Go type would otherwise encode
// it as an empty string.
func (h *CnpgObjectStoreHandler) ToApplicationConfig(component *oam.Component, namespace string) (stack.ApplicationConfig, error) {
	spec, props, err := decodeKindSpec[barmanv1.ObjectStoreSpec](component.Properties, "barmancloud.cnpg.io/v1 ObjectStoreSpec")
	if err != nil {
		return nil, err
	}
	if err := refuseUncarriedSpecValues(props, spec, cnpgDefaultedZeros(cnpgObjectStoreDefaultedZeroFields)); err != nil {
		return nil, err
	}
	cfg := &CnpgObjectStoreConfig{Name: component.Name, ObjectName: componentObjectName(component), Metadata: component.ObjectMetadata(), Namespace: namespace, Spec: *spec}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if err := refuseUnauthoredRequired(props, cnpgObjectStoreRequired); err != nil {
		return nil, err
	}
	return cfg, nil
}

// cnpgObjectStoreRequired is the required list of the cnpg-objectstore kind,
// generated (kind_required.go) as cnpgClusterRequired is: every field the
// ObjectStore CRD requires that the Go type writes whether or not it was
// authored, the name and the key of each Secret reference of the credentials
// among them, and those of the Kubernetes types the sidecar's configuration
// embeds (an environment variable's name, a resource claim's name). Each is
// refused where its parent is authored and it is not.
var cnpgObjectStoreRequired = generatedKindRequired("cnpg-objectstore")

// cnpgObjectStoreRequiredText is what the generated required paths of the
// cnpg-objectstore kind say of themselves (requiredText): the sentence
// validate refuses an empty destination path with, kept byte for byte.
// validate refuses an authored empty one as well, which the generated list
// does not.
var cnpgObjectStoreRequiredText = map[string]string{
	"configuration.destinationPath": cnpgObjectStoreDestinationText,
}

// cnpgObjectStoreDestinationText is what validate's refusal of an empty
// destination path says of it, and what the generated list says of it.
const cnpgObjectStoreDestinationText = "the object store path backups and WAL are written to"

// CnpgObjectStoreConfig implements stack.ApplicationConfig for
// cnpg-objectstore components. Spec is the decoded ObjectStoreSpec exactly as
// authored.
type CnpgObjectStoreConfig struct {
	Name string
	// ObjectName names the ObjectStore (oam.Component.ObjectName). Empty for
	// the application's name.
	ObjectName string
	// Metadata is the labels and annotations authored for the ObjectStore
	// (oam.Component.ObjectMetadata).
	Metadata  oam.ObjectMetadata
	Namespace string
	Spec      barmanv1.ObjectStoreSpec
}

// validate refuses a spec the ObjectStore CRD would refuse for a reason the
// strict decode cannot see: no destination path, or a server name, which the
// shared Barman type carries but the plugin's CRD forbids on an ObjectStore.
func (c *CnpgObjectStoreConfig) validate() error {
	if c.Spec.Configuration.DestinationPath == "" {
		return errors.New("configuration.destinationPath: required (" + cnpgObjectStoreDestinationText + ")")
	}
	if c.Spec.Configuration.ServerName != "" {
		return errors.New("configuration.serverName: not allowed on an ObjectStore (set the serverName plugin parameter in the Cluster that uses it)")
	}
	return nil
}

// ApplyPolicy caps the cpu and memory requests and limits of the plugin
// sidecar, which runs in every instance pod of a Cluster that uses this store,
// at the policy maxima, as cnpg-cluster caps the instance containers. It fills
// no default.
func (c *CnpgObjectStoreConfig) ApplyPolicy(p oam.EnvironmentPolicy) error {
	if p == nil {
		return nil
	}
	if err := enforceMaxContainerResources(c.Spec.InstanceSidecarConfiguration.Resources, p); err != nil {
		return errors.Wrap(err, "instanceSidecarConfiguration.resources")
	}
	return nil
}

// Generate emits the ObjectStore: kure's identity-only constructor plus a deep
// copy of the spec. The parse-time refusals are repeated, since the config is
// exported, and the sidecar's resources get admission's request/limit and
// hugepages checks (validateCnpgResources): the plugin copies them onto a
// container in every instance pod.
func (c *CnpgObjectStoreConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	if err := validateCnpgResources("instanceSidecarConfiguration", c.Spec.InstanceSidecarConfiguration.Resources); err != nil {
		return nil, err
	}
	store := kurecnpg.CreateObjectStore(kindObjectName(c.ObjectName, app.Name), app.Namespace)
	c.Spec.DeepCopyInto(&store.Spec)
	return kindObject(store, c.Metadata)
}
