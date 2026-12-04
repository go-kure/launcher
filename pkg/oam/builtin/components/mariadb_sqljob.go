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

// MariadbSqlJobHandler handles OAM mariadb-sqljob components: the kind-named
// projection of a k8s.mariadb.com/v1alpha1 SqlJob, SQL the mariadb-operator
// runs against a MariaDB as a Job or a CronJob (go-kure/launcher#1819).
//
// Its properties are exactly the top-level fields of mdbv1.SqlJobSpec, under
// their json names, decoded strictly. It emits the SqlJob and nothing else, and
// is held as mariadb-backup is.
type MariadbSqlJobHandler struct{}

// CanHandle returns true for the mariadb-sqljob component type.
func (h *MariadbSqlJobHandler) CanHandle(componentType string) bool {
	return componentType == "mariadb-sqljob"
}

// PropertySchema declares every top-level SqlJobSpec field by its json name, and
// publishes the nested fields the build refuses unauthored (publishNestedRequired).
func (h *MariadbSqlJobHandler) PropertySchema() map[string]oam.PropertySchema {
	return publishNestedRequired("mariadb-sqljob", oam.DeclareBounds(mariadbSchema("SqlJob", mariadbSqlJobProps, mariadbJobNotes),
		mariadbBounds(reflect.TypeFor[mdbv1.SqlJobSpec](), nil)))
}

var mariadbSqlJobKind = &policyHeldKind[mdbv1.SqlJobSpec]{
	policyFreeKind: policyFreeKind[mdbv1.SqlJobSpec]{
		upstream:          "k8s.mariadb.com/v1alpha1 SqlJobSpec",
		generatedRequired: generatedKindRequired("mariadb-sqljob"),
		defaultedZeros:    mariadbJobZeros("backoffLimit", "restartPolicy"),
		build: func(name, namespace string, spec *mdbv1.SqlJobSpec) client.Object {
			obj := &mdbv1.SqlJob{TypeMeta: mariadbTypeMeta("SqlJob"), ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
			spec.DeepCopyInto(&obj.Spec)
			return obj
		},
	},
	enforce: func(spec *mdbv1.SqlJobSpec, p oam.Policy) error { return enforceMariadbWalk(spec, p) },
}

// ToApplicationConfig decodes an OAM mariadb-sqljob component into its config.
func (h *MariadbSqlJobHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return mariadbJobConfig("mariadb-sqljob", mariadbSqlJobKind.config, component)
}

// ContractMetadata declares the mariadb-sqljob kind's contract.
func (h *MariadbSqlJobHandler) ContractMetadata() oam.ContractMetadata {
	return contract("mariadb-sqljob")
}

// ComponentObject declares the mariadb-sqljob kind's SqlJob.
func (h *MariadbSqlJobHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return mariadbKind("SqlJob"), oam.ObjectScopeNamespaced
}

// DeclaredKindScope declares the SqlJob's scope for the object kind check.
func (h *MariadbSqlJobHandler) DeclaredKindScope() (schema.GroupKind, apiextv1.ResourceScope) {
	return mariadbNamespaced("SqlJob")
}
