package components

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	mdbv1 "github.com/mariadb-operator/mariadb-operator/v26/api/v1alpha1"

	"github.com/go-kure/launcher/pkg/oam"
)

// The kind components of the mariadb-operator API (go-kure/launcher#1819) that
// start pods: mariadb, mariadb-backup, mariadb-physicalbackup, mariadb-restore
// and mariadb-sqljob. This file holds what they take from the operator's Go
// types; mariadb_kinds_test.go holds what the environment policy asks of them.

// The linked module and the directory of its CRDs, which the module ships.
const (
	mariadbModulePath = "github.com/mariadb-operator/mariadb-operator/v26"
	mariadbCRDs       = "config/crd/bases/k8s.mariadb.com_"
)

// requiredWrittenWithoutConstructor are the kind components of a CRD-backed API
// whose objects no base-library constructor builds, so that README.md's kind
// inventory, which is the base library's constructors, has no row for them:
// launcher builds the mariadb-operator's objects from the operator's own types.
// TestRequiredWrittenKinds_CoverEveryCRDKind counts them with the inventory's.
var requiredWrittenWithoutConstructor = []string{
	"mariadb", "mariadb-backup", "mariadb-physicalbackup", "mariadb-restore", "mariadb-sqljob",
}

// The defaulted-and-written fields of the job kinds (kind_api_sets_internal_test.go).
var (
	mariadbWaitForItDefault = map[string]string{"mariaDbRef.waitForIt": "true"}
	mariadbSuspendDefault   = map[string]string{"schedule.suspend": "the type writes false, which is the API's own default"}
)

// mariadbBase is the properties a kind builds from: the fields the operator
// requires of it.
func mariadbBase(component string) map[string]any {
	db := map[string]any{"name": "db"}
	switch component {
	case "mariadb":
		return map[string]any{"storage": map[string]any{"size": "1Gi"}}
	case "mariadb-backup", "mariadb-physicalbackup":
		return map[string]any{"mariaDbRef": db, "storage": map[string]any{"volume": map[string]any{"emptyDir": map[string]any{}}}}
	case "mariadb-restore":
		return map[string]any{"mariaDbRef": db, "backupRef": map[string]any{"name": "backup"}}
	}
	return map[string]any{"mariaDbRef": db, "username": "app", "passwordSecretKeyRef": map[string]any{"name": "sql-credentials", "key": "password"}, "sql": "SELECT 1"}
}

// mariadbKinds lists the five kinds with the spec type each decodes into.
var mariadbKinds = []struct {
	component string
	handler   interface {
		PropertySchema() map[string]oam.PropertySchema
	}
	spec  reflect.Type
	props []mariadbProp
}{
	{"mariadb", &MariadbHandler{}, reflect.TypeFor[mdbv1.MariaDBSpec](), mariadbMariaDBProps},
	{"mariadb-backup", &MariadbBackupHandler{}, reflect.TypeFor[mdbv1.BackupSpec](), mariadbBackupProps},
	{"mariadb-physicalbackup", &MariadbPhysicalBackupHandler{}, reflect.TypeFor[mdbv1.PhysicalBackupSpec](), mariadbPhysicalBackupProps},
	{"mariadb-restore", &MariadbRestoreHandler{}, reflect.TypeFor[mdbv1.RestoreSpec](), mariadbRestoreProps},
	{"mariadb-sqljob", &MariadbSqlJobHandler{}, reflect.TypeFor[mdbv1.SqlJobSpec](), mariadbSqlJobProps},
}

// The paths of a MariaDB the generated required list asks for only under an
// authored parent, which the API server accepts left out
// (kindRequiredForced). Each is an optional section whose operator default
// stands in: a Secret the operator generates, an init container image the
// operator chooses.
func init() {
	const generated = "accepted: the operator generates the Secret and its key when the reference is left out"
	const operatorImage = "accepted: the operator runs its own init container image when the section is left out"
	for path, parent := range map[string]string{
		"mariadb galera.agent.basicAuth.passwordSecretKeyRef.key":      "galera.agent.basicAuth.passwordSecretKeyRef",
		"mariadb replication.agent.basicAuth.passwordSecretKeyRef.key": "replication.agent.basicAuth.passwordSecretKeyRef",
		"mariadb metrics.passwordSecretKeyRef.key":                     "metrics.passwordSecretKeyRef",
		"mariadb rootPasswordSecretKeyRef.key":                         "rootPasswordSecretKeyRef",
	} {
		kindRequiredForced[path] = kindForcedParent{parent, generated, nil, false}
	}
	for path, parent := range map[string]string{
		"mariadb galera.initContainer.image":      "galera.initContainer",
		"mariadb replication.initContainer.image": "replication.initContainer",
	} {
		kindRequiredForced[path] = kindForcedParent{parent, operatorImage, nil, false}
	}
}

// mariadbJSONKeys returns the json names of the top-level fields of the spec
// type t, those of an inline struct included, sorted.
func mariadbJSONKeys(t reflect.Type) []string {
	var keys []string
	_ = mariadbFields(t, reflect.Value{}, func(name string, f reflect.StructField, _ reflect.Value) error {
		if name != "" {
			keys = append(keys, name)
			return nil
		}
		keys = append(keys, mariadbJSONKeys(f.Type)...)
		return nil
	})
	slices.Sort(keys)
	return keys
}

// TestMariadbKinds_SchemaCoversSpec: each kind publishes exactly the top-level
// json keys of its operator type, so a field the operator adds, removes or
// renames at a version bump fails here, in either direction, and the table of
// mariadb_schema_table.go is read against the types it describes.
func TestMariadbKinds_SchemaCoversSpec(t *testing.T) {
	for _, k := range mariadbKinds {
		t.Run(k.component, func(t *testing.T) {
			var published []string
			for name := range k.handler.PropertySchema() {
				published = append(published, name)
			}
			slices.Sort(published)
			if want := mariadbJSONKeys(k.spec); !slices.Equal(published, want) {
				t.Errorf("published keys differ from the json tags of %s:\n  published %v\n  type      %v", k.spec.Name(), published, want)
			}
			var table []string
			for _, p := range k.props {
				table = append(table, p.name)
			}
			slices.Sort(table)
			if !slices.Equal(table, published) {
				t.Errorf("the table of mariadb_schema_table.go lists %v, not the published keys %v", table, published)
			}
		})
	}
}

// TestMariadbKinds_WalkPlaces pins the places the policy walk reaches, per
// kind, each with the classes it can raise. A new place that a dependency bump
// brings (a nested object with its own resources, a claim, a host path) shows
// as a failing line here: read it, and add it to the list when the policy
// should hold it, which it does by default, since the walk is by type.
func TestMariadbKinds_WalkPlaces(t *testing.T) {
	want := map[string][]string{
		"mariadb": {
			"bootstrapFrom.restoreJob.resources: resource-maximum",
			"bootstrapFrom.stagingStorage.persistentVolumeClaim: storage-maximum",
			"bootstrapFrom.stagingStorage.volume.hostPath: host-path",
			"bootstrapFrom.volume.hostPath: host-path",
			"galera.agent.resources: resource-maximum",
			"galera.agent.securityContext: container-capability,privileged",
			"galera.config.volumeClaimTemplate: storage-maximum",
			"galera.initContainer.resources: resource-maximum",
			"galera.initContainer.securityContext: container-capability,privileged",
			"galera.initJob.resources: resource-maximum",
			"galera.recovery.job.resources: resource-maximum",
			"initContainers[].resources: resource-maximum",
			"metrics.exporter.resources: resource-maximum",
			"metrics.exporter.securityContext: container-capability,privileged",
			"replication.agent.resources: resource-maximum",
			"replication.agent.securityContext: container-capability,privileged",
			"replication.initContainer.resources: resource-maximum",
			"replication.initContainer.securityContext: container-capability,privileged",
			"replication.replica.bootstrapFrom.restoreJob.resources: resource-maximum",
			"resources: resource-maximum",
			"securityContext: container-capability,privileged",
			"sidecarContainers[].resources: resource-maximum",
			"storage: storage-maximum",
			"storage.volumeClaimTemplate: storage-maximum",
			"volumes[].ephemeral.volumeClaimTemplate: storage-maximum",
			"volumes[].hostPath: host-path",
		},
		"mariadb-backup": {
			"resources: resource-maximum",
			"securityContext: container-capability,privileged",
			"stagingStorage.persistentVolumeClaim: storage-maximum",
			"stagingStorage.volume.hostPath: host-path",
			"storage.persistentVolumeClaim: storage-maximum",
			"storage.volume.hostPath: host-path",
		},
	}
	want["mariadb-physicalbackup"] = want["mariadb-backup"]
	want["mariadb-restore"] = []string{
		"resources: resource-maximum",
		"securityContext: container-capability,privileged",
		"stagingStorage.persistentVolumeClaim: storage-maximum",
		"stagingStorage.volume.hostPath: host-path",
		"volume.hostPath: host-path",
	}
	want["mariadb-sqljob"] = []string{
		"resources: resource-maximum",
		"securityContext: container-capability,privileged",
	}
	for _, k := range mariadbKinds {
		t.Run(k.component, func(t *testing.T) {
			got := mariadbWalkPlaces(k.spec)
			if !slices.Equal(got, want[k.component]) {
				t.Errorf("places of %s:\n  got  %s\n  want %s", k.spec.Name(), strings.Join(got, "\n       "), strings.Join(want[k.component], "\n       "))
			}
		})
	}
}

// TestMariadbKinds_BoundsAreTheWalks: a class is declared on a top-level
// property exactly where the walk, or the image and replica checks, can raise
// it, so the schema never declares a bound the build cannot refuse nor leaves
// a refusal undeclared.
func TestMariadbKinds_BoundsAreTheWalks(t *testing.T) {
	declared := func(props map[string]oam.PropertySchema) map[string][]oam.RefusalClass {
		out := map[string][]oam.RefusalClass{}
		for name, p := range props {
			if len(p.BoundedBy) > 0 {
				out[name] = slices.Clone(p.BoundedBy)
			}
		}
		return out
	}
	want := mariadbBounds(reflect.TypeFor[mdbv1.MariaDBSpec](), mariadbBoundsExtra)
	got := declared((&MariadbHandler{}).PropertySchema())
	for name, classes := range want {
		if !slices.Equal(slices.Sorted(slices.Values(got[name])), slices.Sorted(slices.Values(classes))) {
			t.Errorf("mariadb %s: declared %v, want %v", name, got[name], classes)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("mariadb %s declares %v, which nothing raises", name, got[name])
		}
	}
	for _, name := range []string{"image", "replicas", "storage", "volumes", "resources", "securityContext", "initContainers", "sidecarContainers", "metrics", "galera", "replication", "bootstrapFrom"} {
		if len(got[name]) == 0 {
			t.Errorf("mariadb %s declares no bound", name)
		}
	}
}
