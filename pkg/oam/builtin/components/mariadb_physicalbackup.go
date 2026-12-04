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

// MariadbPhysicalBackupHandler handles OAM mariadb-physicalbackup components:
// the kind-named projection of a k8s.mariadb.com/v1alpha1 PhysicalBackup, a
// physical (file level) backup the mariadb-operator runs as a Job, a CronJob or
// a volume snapshot (go-kure/launcher#1819).
//
// Its properties are exactly the top-level fields of mdbv1.PhysicalBackupSpec,
// under their json names, decoded strictly. It emits the PhysicalBackup and
// nothing else, and is held as mariadb-backup is.
type MariadbPhysicalBackupHandler struct{}

// CanHandle returns true for the mariadb-physicalbackup component type.
func (h *MariadbPhysicalBackupHandler) CanHandle(componentType string) bool {
	return componentType == "mariadb-physicalbackup"
}

// PropertySchema declares every top-level PhysicalBackupSpec field by its json
// name, and publishes the nested fields the build refuses unauthored
// (publishNestedRequired).
func (h *MariadbPhysicalBackupHandler) PropertySchema() map[string]oam.PropertySchema {
	return publishNestedRequired("mariadb-physicalbackup", oam.DeclareBounds(mariadbSchema("PhysicalBackup", mariadbPhysicalBackupProps, mariadbJobNotes),
		mariadbBounds(reflect.TypeFor[mdbv1.PhysicalBackupSpec](), nil)))
}

var mariadbPhysicalBackupKind = &policyHeldKind[mdbv1.PhysicalBackupSpec]{
	policyFreeKind: policyFreeKind[mdbv1.PhysicalBackupSpec]{
		upstream:          "k8s.mariadb.com/v1alpha1 PhysicalBackupSpec",
		generatedRequired: generatedKindRequired("mariadb-physicalbackup"),
		// The operator skips the rest of its defaults, backoffLimit and
		// compression included, for a backup of volume snapshots
		// (PhysicalBackup.SetDefaults in operator 26.10.2), so a zero there
		// changes nothing; the CRD's defaults apply to both.
		defaultedZerosFor: func(spec *mdbv1.PhysicalBackupSpec) defaultedZeroFields {
			if spec.Storage.VolumeSnapshot != nil {
				return mariadbJobZeros("restartPolicy", "logLevel")
			}
			return mariadbJobZeros("backoffLimit", "restartPolicy", "logLevel", "compression")
		},
		build: func(name, namespace string, spec *mdbv1.PhysicalBackupSpec) client.Object {
			obj := &mdbv1.PhysicalBackup{TypeMeta: mariadbTypeMeta("PhysicalBackup"), ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
			spec.DeepCopyInto(&obj.Spec)
			return obj
		},
	},
	enforce: func(spec *mdbv1.PhysicalBackupSpec, p oam.Policy) error { return enforceMariadbWalk(spec, p) },
}

// ToApplicationConfig decodes an OAM mariadb-physicalbackup component into its config.
func (h *MariadbPhysicalBackupHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return mariadbJobConfig("mariadb-physicalbackup", mariadbPhysicalBackupKind.config, component)
}

// ContractMetadata declares the mariadb-physicalbackup kind's contract.
func (h *MariadbPhysicalBackupHandler) ContractMetadata() oam.ContractMetadata {
	return contract("mariadb-physicalbackup")
}

// ComponentObject declares the mariadb-physicalbackup kind's PhysicalBackup.
func (h *MariadbPhysicalBackupHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return mariadbKind("PhysicalBackup"), oam.ObjectScopeNamespaced
}

// DeclaredKindScope declares the PhysicalBackup's scope for the object kind check.
func (h *MariadbPhysicalBackupHandler) DeclaredKindScope() (schema.GroupKind, apiextv1.ResourceScope) {
	return mariadbNamespaced("PhysicalBackup")
}
