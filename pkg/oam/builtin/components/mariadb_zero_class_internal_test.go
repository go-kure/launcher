package components

import (
	"encoding/json"
	"slices"
	"testing"

	mdbv1 "github.com/mariadb-operator/mariadb-operator/v26/api/v1alpha1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
)

// The class of the defaulted zero (go-kure/launcher#1826): a scalar the author
// writes as 0, "" or false that the operator's type omits, or that the
// operator's SetDefaults reads as unset, so a default takes its place. These
// tests hold the five kinds' lists against both sources of such a default:
// every non-zero default of the kind's CRD, read mechanically, and the fields the
// operator's own SetDefaults fills over a zero, swept by hand from the pinned
// module and listed here.

// mariadbZeroListsOf is, for each kind, the keys of the largest list the kind
// refuses: every conditional section enabled, no volume snapshots.
func mariadbZeroListsOf() map[string][]string {
	keys := func(z defaultedZeroFields) []string {
		var out []string
		for k := range z.fields {
			out = append(out, k)
		}
		slices.Sort(out)
		return out
	}
	all := &mdbv1.MariaDBSpec{
		BootstrapFrom: &mdbv1.BootstrapFrom{},
		Metrics:       &mdbv1.MariadbMetrics{Enabled: true},
		Galera:        &mdbv1.Galera{Enabled: true, GaleraSpec: mdbv1.GaleraSpec{Agent: mdbv1.Agent{BasicAuth: &mdbv1.BasicAuth{Enabled: true}}}},
		Replication:   &mdbv1.Replication{Enabled: true, ReplicationSpec: mdbv1.ReplicationSpec{Agent: mdbv1.Agent{BasicAuth: &mdbv1.BasicAuth{Enabled: true}}}},
	}
	return map[string][]string{
		"mariadb":                keys(mariadbZerosOf(all)),
		"mariadb-backup":         keys(mariadbBackupKind.defaultedZeros),
		"mariadb-physicalbackup": keys(mariadbPhysicalBackupKind.defaultedZerosFor(&mdbv1.PhysicalBackupSpec{})),
		"mariadb-restore":        keys(mariadbRestoreKind.defaultedZeros),
		"mariadb-sqljob":         keys(mariadbSqlJobKind.defaultedZeros),
	}
}

// crdNonZeroDefaults lists the path (from the spec, [] into an array) of each
// scalar of a CRD schema whose default is neither 0, false nor "".
func crdNonZeroDefaults(s apiextensionsv1.JSONSchemaProps, at string, out *[]string) {
	if s.Default != nil {
		var v any
		if err := json.Unmarshal(s.Default.Raw, &v); err == nil {
			switch d := v.(type) {
			case string:
				if d != "" {
					*out = append(*out, at)
				}
			case float64:
				if d != 0 {
					*out = append(*out, at)
				}
			case bool:
				if d {
					*out = append(*out, at)
				}
			}
		}
	}
	for name, p := range s.Properties {
		child := name
		if at != "" {
			child = at + "." + name
		}
		crdNonZeroDefaults(p, child, out)
	}
	if s.Items != nil && s.Items.Schema != nil {
		crdNonZeroDefaults(*s.Items.Schema, at+"[]", out)
	}
}

// mariadbCRDDefaultsHandledElsewhere are the CRD defaults a list does not hold.
var mariadbCRDDefaultsHandledElsewhere = map[string]string{
	"mariaDbRef.waitForIt": "the job kinds fill it before the decode (withMariadbRefDefault)",
}

// TestMariadbKinds_EveryCRDDefaultIsHeld: each non-zero default of a kind's CRD
// is on its defaulted-zero list, or named as handled elsewhere. A default a
// module bump adds fails here until it is classified.
func TestMariadbKinds_EveryCRDDefaultIsHeld(t *testing.T) {
	lists := mariadbZeroListsOf()
	for kind, list := range lists {
		crd := generatedKindCRDOf(t, kind)
		if crd == nil {
			t.Fatalf("no CRD for %s", kind)
		}
		spec := crd.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"]
		var defaults []string
		crdNonZeroDefaults(spec, "", &defaults)
		if len(defaults) == 0 {
			t.Fatalf("%s: the CRD walk found no default at all: the control failed", kind)
		}
		for _, path := range defaults {
			if _, ok := mariadbCRDDefaultsHandledElsewhere[path]; ok {
				continue
			}
			if !slices.Contains(list, path) {
				t.Errorf("%s: the CRD defaults %s to a non-zero value and the kind's defaulted-zero list does not hold it (list: %v)", kind, path, list)
			}
		}
	}
}

// mariadbOperatorFills are the fields the operator's SetDefaults chain fills
// over a zero, empty or unset scalar of each kind, swept by hand from
// api/v1alpha1 of operator 26.10.2 (MariaDB.SetDefaults, Galera, Replication and
// Agent, BasicAuth, BootstrapFrom, UpdateStrategy; Backup, PhysicalBackup,
// Restore and SqlJob SetDefaults). A pointer field is no member: a zero behind a
// pointer is carried, and the default fills only a nil.
// "refused by" says where the kind refuses it when its list does not.
var mariadbOperatorFills = map[string]map[string]string{
	"mariadb": {
		"port": "", "replicas": "", "metrics.exporter.port": "", "metrics.username": "",
		"image": "", "metrics.exporter.image": "", "galera.agent.image": "",
		"replication.agent.image": "",
		"galera.agent.port":       "", "galera.agent.probePort": "", "galera.agent.basicAuth.username": "",
		"galera.replicaThreads": "", "galera.sst": "", "galera.galeraLibPath": "",
		"replication.agent.port": "", "replication.agent.probePort": "", "replication.agent.basicAuth.username": "",
		"bootstrapFrom.backupContentType": "", "updateStrategy.type": "",
	},
	"mariadb-backup":         {"backoffLimit": "", "compression": "", "maxRetention": "refuseZeroMaxRetention"},
	"mariadb-physicalbackup": {"backoffLimit": "", "compression": "", "maxRetention": "refuseZeroMaxRetention"},
	"mariadb-restore":        {"backoffLimit": ""},
	"mariadb-sqljob":         {"backoffLimit": ""},
}

// TestMariadbKinds_EveryOperatorFillIsHeld: each field the operator's own
// SetDefaults fills over a zero is on the kind's list or refused where the table
// says.
func TestMariadbKinds_EveryOperatorFillIsHeld(t *testing.T) {
	lists := mariadbZeroListsOf()
	for kind, fills := range mariadbOperatorFills {
		for path, by := range fills {
			if by != "" {
				continue
			}
			if !slices.Contains(lists[kind], path) {
				t.Errorf("%s: the operator fills %s over a zero or empty value and the kind's defaulted-zero list does not hold it (list: %v)", kind, path, lists[kind])
			}
		}
	}
}
