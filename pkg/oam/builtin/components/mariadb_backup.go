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

// MariadbBackupHandler handles OAM mariadb-backup components: the kind-named
// projection of a k8s.mariadb.com/v1alpha1 Backup, a logical backup the
// mariadb-operator runs as a Job (or a CronJob, with `schedule`)
// (go-kure/launcher#1819).
//
// Its properties are exactly the top-level fields of mdbv1.BackupSpec, under
// their json names, decoded strictly. It emits the Backup and nothing else.
// The Job's pod is held by the walk in mariadb_common.go: its cpu and memory,
// its security context, the storage request of a claim it names and a host
// path volume. It names no image: the job pods run the image of the MariaDB the
// Backup refers to and also the operator's own image, chosen in the operator's
// configuration; launcher's registry policy does not see either.
type MariadbBackupHandler struct{}

// CanHandle returns true for the mariadb-backup component type.
func (h *MariadbBackupHandler) CanHandle(componentType string) bool {
	return componentType == "mariadb-backup"
}

// PropertySchema declares every top-level BackupSpec field by its json name, and
// publishes the nested fields the build refuses unauthored (publishNestedRequired).
func (h *MariadbBackupHandler) PropertySchema() map[string]oam.PropertySchema {
	return publishNestedRequired("mariadb-backup", oam.DeclareBounds(mariadbSchema("Backup", mariadbBackupProps, mariadbJobNotes),
		mariadbBounds(reflect.TypeFor[mdbv1.BackupSpec](), nil)))
}

var mariadbBackupKind = &policyHeldKind[mdbv1.BackupSpec]{
	policyFreeKind: policyFreeKind[mdbv1.BackupSpec]{
		upstream:          "k8s.mariadb.com/v1alpha1 BackupSpec",
		generatedRequired: generatedKindRequired("mariadb-backup"),
		defaultedZeros:    mariadbJobZeros("backoffLimit", "restartPolicy", "logLevel", "compression"),
		build: func(name, namespace string, spec *mdbv1.BackupSpec) client.Object {
			obj := &mdbv1.Backup{TypeMeta: mariadbTypeMeta("Backup"), ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
			spec.DeepCopyInto(&obj.Spec)
			return obj
		},
	},
	enforce: func(spec *mdbv1.BackupSpec, p oam.Policy) error { return enforceMariadbWalk(spec, p) },
}

// ToApplicationConfig decodes an OAM mariadb-backup component into its config.
func (h *MariadbBackupHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return mariadbJobConfig("mariadb-backup", mariadbBackupKind.config, component)
}

// ContractMetadata declares the mariadb-backup kind's contract.
func (h *MariadbBackupHandler) ContractMetadata() oam.ContractMetadata {
	return contract("mariadb-backup")
}

// ComponentObject declares the mariadb-backup kind's Backup.
func (h *MariadbBackupHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return mariadbKind("Backup"), oam.ObjectScopeNamespaced
}

// DeclaredKindScope declares the Backup's scope for the object kind check.
func (h *MariadbBackupHandler) DeclaredKindScope() (schema.GroupKind, apiextv1.ResourceScope) {
	return mariadbNamespaced("Backup")
}
