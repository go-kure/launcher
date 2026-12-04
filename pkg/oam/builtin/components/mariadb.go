package components

import (
	"reflect"

	"github.com/go-kure/kure/pkg/stack"
	mdbv1 "github.com/mariadb-operator/mariadb-operator/v26/api/v1alpha1"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
)

// MariadbHandler handles OAM mariadb components: the kind-named projection of
// a k8s.mariadb.com/v1alpha1 MariaDB, the database server the mariadb-operator
// runs as a StatefulSet (go-kure/launcher#1819).
//
// Its properties are exactly the top-level fields of mdbv1.MariaDBSpec, under
// their json names, decoded strictly (decodeKindSpec). It emits the MariaDB,
// named after the component unless `objectName` names it, in the build
// namespace, and nothing else. The environment policy holds the instance count,
// the image of every container the operator starts for it, and every place of
// the walk in mariadb_common.go.
type MariadbHandler struct{}

// CanHandle returns true for the mariadb component type.
func (h *MariadbHandler) CanHandle(componentType string) bool {
	return componentType == "mariadb"
}

// mariadbBoundsExtra are the classes of the properties that name an image or
// the instance count, which the walk does not reach: it reads types, and these
// are plain strings and numbers.
var mariadbBoundsExtra = map[string][]oam.RefusalClass{
	"replicas":       {oam.RefusalReplicaMaximum},
	"image":          {oam.RefusalRegistry},
	"initContainers": {oam.RefusalRegistry},
	// The images of the exporter and of the agent and init container of
	// replication and galera sit below these three.
	"metrics":           {oam.RefusalRegistry},
	"replication":       {oam.RefusalRegistry},
	"galera":            {oam.RefusalRegistry},
	"sidecarContainers": {oam.RefusalRegistry},
}

// PropertySchema declares every top-level MariaDBSpec field by its json name, and
// publishes the nested fields the build refuses unauthored (publishNestedRequired).
func (h *MariadbHandler) PropertySchema() map[string]oam.PropertySchema {
	notes := map[string]string{
		"replicas": "Held to the policy's replica maximum.",
		"image":    "Under a registry allowlist it is held to it, and an image left out is refused, since the operator then chooses the image.",
		"storage":  "Its size and the storage request of its volumeClaimTemplate are held to the policy's storage maximum.",
		"volumes":  "A hostPath volume is refused unless the policy allows host paths; the storage request of an ephemeral volume's claim is held to the storage maximum.",
	}
	return publishNestedRequired("mariadb", oam.DeclareBounds(
		mariadbSchema("MariaDB", mariadbMariaDBProps, notes),
		mariadbBounds(reflect.TypeFor[mdbv1.MariaDBSpec](), mariadbBoundsExtra)))
}

// mariadbKindValue is the mariadb kind: see policyHeldKind. The CRD requires no
// field at the top level of the spec, so a document with no `storage` builds
// with `storage: {}`, which the operator then defaults; the fields the CRD
// requires below an authored section are held by the generated required list.
var mariadbKindValue = &policyHeldKind[mdbv1.MariaDBSpec]{
	policyFreeKind: policyFreeKind[mdbv1.MariaDBSpec]{
		upstream:          "k8s.mariadb.com/v1alpha1 MariaDBSpec",
		generatedRequired: generatedKindRequired("mariadb"),
		defaultedZerosFor: mariadbZerosOf,
		validate: func(spec *mdbv1.MariaDBSpec) error {
			return validateMariadbImages(spec, oam.ImageLevelTagged)
		},
		validateAt: validateMariadbImages,
		images:     mariadbImageReferences,
		build: func(name, namespace string, spec *mdbv1.MariaDBSpec) client.Object {
			obj := &mdbv1.MariaDB{TypeMeta: mariadbTypeMeta("MariaDB"), ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
			spec.DeepCopyInto(&obj.Spec)
			return obj
		},
	},
	enforce: enforceMariadb,
}

// ToApplicationConfig decodes an OAM mariadb component into its config. The
// object takes the namespace of the application it is generated in.
func (h *MariadbHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	if err := refuseEmptyInitContainerImages(component); err != nil {
		return nil, err
	}
	return mariadbKindValue.config(component)
}

// ContractMetadata declares the mariadb kind's contract.
func (h *MariadbHandler) ContractMetadata() oam.ContractMetadata { return contract("mariadb") }

// ComponentObject declares the mariadb kind's MariaDB.
func (h *MariadbHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return mariadbKind("MariaDB"), oam.ObjectScopeNamespaced
}

// DeclaredKindScope declares the MariaDB's scope for the object kind check.
func (h *MariadbHandler) DeclaredKindScope() (schema.GroupKind, apiextv1.ResourceScope) {
	return mariadbNamespaced("MariaDB")
}
