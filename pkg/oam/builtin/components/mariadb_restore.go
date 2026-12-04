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

// MariadbRestoreHandler handles OAM mariadb-restore components: the kind-named
// projection of a k8s.mariadb.com/v1alpha1 Restore, a restore the
// mariadb-operator runs as a Job (go-kure/launcher#1819).
//
// Its properties are exactly the top-level fields of mdbv1.RestoreSpec, under
// their json names, decoded strictly. It emits the Restore and nothing else,
// and is held as mariadb-backup is.
type MariadbRestoreHandler struct{}

// CanHandle returns true for the mariadb-restore component type.
func (h *MariadbRestoreHandler) CanHandle(componentType string) bool {
	return componentType == "mariadb-restore"
}

// PropertySchema declares every top-level RestoreSpec field by its json name, and
// publishes the nested fields the build refuses unauthored (publishNestedRequired).
func (h *MariadbRestoreHandler) PropertySchema() map[string]oam.PropertySchema {
	return publishNestedRequired("mariadb-restore", oam.DeclareBounds(mariadbSchema("Restore", mariadbRestoreProps, mariadbJobNotes),
		mariadbBounds(reflect.TypeFor[mdbv1.RestoreSpec](), nil)))
}

var mariadbRestoreKind = &policyHeldKind[mdbv1.RestoreSpec]{
	policyFreeKind: policyFreeKind[mdbv1.RestoreSpec]{
		upstream:          "k8s.mariadb.com/v1alpha1 RestoreSpec",
		generatedRequired: generatedKindRequired("mariadb-restore"),
		defaultedZeros:    mariadbJobZeros("backoffLimit", "restartPolicy", "logLevel"),
		build: func(name, namespace string, spec *mdbv1.RestoreSpec) client.Object {
			obj := &mdbv1.Restore{TypeMeta: mariadbTypeMeta("Restore"), ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
			spec.DeepCopyInto(&obj.Spec)
			return obj
		},
	},
	enforce: func(spec *mdbv1.RestoreSpec, p oam.Policy) error { return enforceMariadbWalk(spec, p) },
}

// ToApplicationConfig decodes an OAM mariadb-restore component into its config.
func (h *MariadbRestoreHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return mariadbJobConfig("mariadb-restore", mariadbRestoreKind.config, component)
}

// ContractMetadata declares the mariadb-restore kind's contract.
func (h *MariadbRestoreHandler) ContractMetadata() oam.ContractMetadata {
	return contract("mariadb-restore")
}

// ComponentObject declares the mariadb-restore kind's Restore.
func (h *MariadbRestoreHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return mariadbKind("Restore"), oam.ObjectScopeNamespaced
}

// DeclaredKindScope declares the Restore's scope for the object kind check.
func (h *MariadbRestoreHandler) DeclaredKindScope() (schema.GroupKind, apiextv1.ResourceScope) {
	return mariadbNamespaced("Restore")
}
